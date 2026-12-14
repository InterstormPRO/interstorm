package dto

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// --- forms -----------------------------------------------------------------

// DocautoFormResponse is one form of the builder. Fields and rules are the
// editable draft; a block only ever runs a published version of them.
type DocautoFormResponse struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	OutputFormat string     `json:"output_format"`
	Status       string     `json:"status"`
	ParentFormID *uuid.UUID `json:"parent_form_id,omitempty"`
	// TemplateFileID is the marked-up template the filler writes into;
	// SourceFileID is the original upload the editor can reset back to.
	TemplateFileID    *uuid.UUID          `json:"template_file_id,omitempty"`
	SourceFileID      *uuid.UUID          `json:"source_file_id,omitempty"`
	Fields            []docautodom.Field  `json:"fields"`
	Repeats           []docautodom.Repeat `json:"repeats"`
	Rules             []docautodom.Rule   `json:"rules"`
	CoverageThreshold int                 `json:"coverage_threshold"`
	// JSONTemplate is the uploaded JSON structure a json form's output
	// repeats, as the user uploaded it (key order is the output's order).
	JSONTemplate json.RawMessage `json:"json_template,omitempty"`
	CreatedBy    *uuid.UUID      `json:"created_by,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

// DocautoFormFromEntity projects a form onto its API shape.
func DocautoFormFromEntity(f *docautodom.Form) DocautoFormResponse {
	fields := f.Fields
	if fields == nil {
		fields = []docautodom.Field{}
	}
	rules := f.Rules
	if rules == nil {
		rules = []docautodom.Rule{}
	}
	repeats := f.Repeats
	if repeats == nil {
		repeats = []docautodom.Repeat{}
	}
	return DocautoFormResponse{
		ID:                f.ID,
		Name:              f.Name,
		Description:       f.Description,
		OutputFormat:      string(f.OutputFormat),
		Status:            string(f.Status),
		ParentFormID:      f.ParentFormID,
		TemplateFileID:    f.TemplateFileID,
		SourceFileID:      f.SourceFileID,
		Fields:            fields,
		Repeats:           repeats,
		Rules:             rules,
		CoverageThreshold: f.CoverageThreshold,
		JSONTemplate:      f.JSONTemplate,
		CreatedBy:         f.CreatedBy,
		CreatedAt:         f.CreatedAt,
		UpdatedAt:         f.UpdatedAt,
	}
}

// DocautoFormsFromEntities projects a list of forms.
func DocautoFormsFromEntities(forms []*docautodom.Form) []DocautoFormResponse {
	out := make([]DocautoFormResponse, 0, len(forms))
	for _, f := range forms {
		out = append(out, DocautoFormFromEntity(f))
	}
	return out
}

// DocautoFormVersionResponse is one immutable published version.
// MissingTemplateTokens lists the field placeholders the template does not
// contain; it is only set on the publish response, where the editor shows it
// as a warning.
type DocautoFormVersionResponse struct {
	ID                    uuid.UUID          `json:"id"`
	FormID                uuid.UUID          `json:"form_id"`
	Version               int                `json:"version"`
	OutputFormat          string             `json:"output_format"`
	TemplateFileID        *uuid.UUID         `json:"template_file_id,omitempty"`
	Fields                []docautodom.Field `json:"fields"`
	Rules                 []docautodom.Rule  `json:"rules"`
	PublishedBy           *uuid.UUID         `json:"published_by,omitempty"`
	PublishedAt           time.Time          `json:"published_at"`
	MissingTemplateTokens []string           `json:"missing_template_tokens,omitempty"`
}

// DocautoFormVersionFromEntity projects a published version.
func DocautoFormVersionFromEntity(v *docautodom.FormVersion) DocautoFormVersionResponse {
	return DocautoFormVersionResponse{
		ID:             v.ID,
		FormID:         v.FormID,
		Version:        v.Version,
		OutputFormat:   string(v.OutputFormat),
		TemplateFileID: v.TemplateFileID,
		Fields:         v.Fields,
		Rules:          v.Rules,
		PublishedBy:    v.PublishedBy,
		PublishedAt:    v.PublishedAt,
	}
}

// DocautoTemplateUpload carries the file part of a multipart form request.
// It is empty for a JSON request.
type DocautoTemplateUpload struct {
	FileName    string
	ContentType string
	Data        []byte
}

// CreateDocautoFormRequest is the draft a user (or an agent through MCP)
// submits. A docx/xlsx form needs the template in the same request; a JSON
// form needs only the field mapping and, optionally, the JSON structure its
// output has to repeat.
type CreateDocautoFormRequest struct {
	Name              string              `json:"name"`
	Description       string              `json:"description"`
	OutputFormat      string              `json:"output_format"`
	ParentFormID      *uuid.UUID          `json:"parent_form_id"`
	Fields            []docautodom.Field  `json:"fields"`
	Repeats           []docautodom.Repeat `json:"repeats"`
	Rules             []docautodom.Rule   `json:"rules"`
	CoverageThreshold int                 `json:"coverage_threshold"`
	JSONTemplate      json.RawMessage     `json:"json_template"`
}

// ToInput combines the JSON body with the uploaded template.
func (r CreateDocautoFormRequest) ToInput(tpl DocautoTemplateUpload) docautodom.FormInput {
	return docautodom.FormInput{
		Name:                r.Name,
		Description:         r.Description,
		OutputFormat:        docautodom.OutputFormat(r.OutputFormat),
		ParentFormID:        r.ParentFormID,
		Fields:              r.Fields,
		Repeats:             r.Repeats,
		Rules:               r.Rules,
		CoverageThreshold:   r.CoverageThreshold,
		TemplateFileName:    tpl.FileName,
		TemplateContentType: tpl.ContentType,
		Template:            tpl.Data,
		JSONTemplate:        r.JSONTemplate,
	}
}

// UpdateDocautoFormRequest patches the draft. Nil members stay untouched, so
// renaming a form does not have to resend its whole field list.
type UpdateDocautoFormRequest struct {
	Name              *string              `json:"name"`
	Description       *string              `json:"description"`
	Fields            *[]docautodom.Field  `json:"fields"`
	Repeats           *[]docautodom.Repeat `json:"repeats"`
	Rules             *[]docautodom.Rule   `json:"rules"`
	CoverageThreshold *int                 `json:"coverage_threshold"`
	JSONTemplate      json.RawMessage      `json:"json_template"`
	ClearJSONTemplate bool                 `json:"clear_json_template"`
	ClearTemplate     bool                 `json:"clear_template"`
}

// ToInput combines the patch with the uploaded template.
func (r UpdateDocautoFormRequest) ToInput(tpl DocautoTemplateUpload) docautodom.FormDraftInput {
	return docautodom.FormDraftInput{
		Name:                r.Name,
		Description:         r.Description,
		Fields:              r.Fields,
		Repeats:             r.Repeats,
		Rules:               r.Rules,
		CoverageThreshold:   r.CoverageThreshold,
		TemplateFileName:    tpl.FileName,
		TemplateContentType: tpl.ContentType,
		Template:            tpl.Data,
		ClearTemplate:       r.ClearTemplate,
		JSONTemplate:        r.JSONTemplate,
		ClearJSONTemplate:   r.ClearJSONTemplate,
	}
}

// --- markup (Studio) -------------------------------------------------------

// DocautoMarkupResponse is the editor's view of a template: every addressable
// block in body order, the fields it can place, and whether the canvas has a
// rendered page to draw on.
type DocautoMarkupResponse struct {
	OutputFormat string                   `json:"output_format"`
	Blocks       []docautodom.MarkupBlock `json:"blocks"`
	Fields       []docautodom.Field       `json:"fields"`
	Repeats      []docautodom.Repeat      `json:"repeats"`
	Preview      bool                     `json:"preview"`
	Aligned      bool                     `json:"aligned"`
}

// DocautoMarkupFromEntity projects a markup map.
func DocautoMarkupFromEntity(m *docautodom.MarkupMap) DocautoMarkupResponse {
	blocks := m.Blocks
	if blocks == nil {
		blocks = []docautodom.MarkupBlock{}
	}
	fields := m.Fields
	if fields == nil {
		fields = []docautodom.Field{}
	}
	repeats := m.Repeats
	if repeats == nil {
		repeats = []docautodom.Repeat{}
	}
	return DocautoMarkupResponse{
		OutputFormat: string(m.Format),
		Blocks:       blocks,
		Fields:       fields,
		Repeats:      repeats,
		Preview:      m.Preview,
		Aligned:      m.Aligned,
	}
}

// DocautoMarkFieldRequest places a field's placeholder over a selection.
// Offset and Length are rune positions in the block's text, which is what the
// browser's selection gives.
type DocautoMarkFieldRequest struct {
	FieldKey string `json:"field_key"`
	BlockID  string `json:"block_id"`
	Offset   int    `json:"offset"`
	Length   int    `json:"length"`
}

// ToEdit converts the request into a domain edit.
func (r DocautoMarkFieldRequest) ToEdit() docautodom.MarkupTokenEdit {
	return docautodom.MarkupTokenEdit{
		FieldKey: r.FieldKey,
		BlockID:  r.BlockID,
		Offset:   r.Offset,
		Length:   r.Length,
	}
}

// DocautoBindPathRequest points a json form's field at a JSON template path.
type DocautoBindPathRequest struct {
	FieldKey string `json:"field_key"`
	Path     string `json:"path"`
}

// ToBinding converts the request into a domain binding.
func (r DocautoBindPathRequest) ToBinding() docautodom.MarkupJSONBinding {
	return docautodom.MarkupJSONBinding{FieldKey: r.FieldKey, Path: r.Path}
}

// DocautoMarkRepeatRequest turns a template row into a repeating group. Group
// is created in the draft when it does not exist yet.
type DocautoMarkRepeatRequest struct {
	Group   string `json:"group"`
	BlockID string `json:"block_id"`
}

// ToEdit converts the request into a domain edit.
func (r DocautoMarkRepeatRequest) ToEdit() docautodom.MarkupRepeatEdit {
	return docautodom.MarkupRepeatEdit{Group: r.Group, BlockID: r.BlockID}
}

// DocautoMarkupSuggestionResponse is one place in the template the system
// worked out for a field. Reason and Confidence say which rule fired and how
// much the user should trust it before applying; Snippet is the template text
// the guess points at, which is what makes the guess checkable.
type DocautoMarkupSuggestionResponse struct {
	FieldKey   string `json:"field_key"`
	BlockID    string `json:"block_id,omitempty"`
	Path       string `json:"path,omitempty"`
	Offset     int    `json:"offset"`
	Length     int    `json:"length"`
	Snippet    string `json:"snippet,omitempty"`
	Reason     string `json:"reason"`
	Confidence int    `json:"confidence"`
	Repeat     string `json:"repeat,omitempty"`
	RepeatRow  string `json:"repeat_row,omitempty"`
}

// DocautoMarkupSuggestionsResponse is the preview of an automatic markup:
// what was found, what was already marked and what was left for a human or a
// model. The three together are the honest "7 of 11" the editor shows.
type DocautoMarkupSuggestionsResponse struct {
	Suggestions []DocautoMarkupSuggestionResponse `json:"suggestions"`
	Placed      []string                          `json:"placed"`
	Unresolved  []string                          `json:"unresolved"`
}

// DocautoMarkupSuggestionsFromEntity projects the matcher's result. The lists
// are never nil: the editor reads them as arrays.
func DocautoMarkupSuggestionsFromEntity(s *docautodom.MarkupSuggestions) DocautoMarkupSuggestionsResponse {
	out := DocautoMarkupSuggestionsResponse{
		Suggestions: make([]DocautoMarkupSuggestionResponse, 0, len(s.Suggestions)),
		Placed:      s.Placed,
		Unresolved:  s.Unresolved,
	}
	if out.Placed == nil {
		out.Placed = []string{}
	}
	if out.Unresolved == nil {
		out.Unresolved = []string{}
	}
	for _, suggestion := range s.Suggestions {
		out.Suggestions = append(out.Suggestions, DocautoMarkupSuggestionResponse{
			FieldKey:   suggestion.FieldKey,
			BlockID:    suggestion.BlockID,
			Path:       suggestion.Path,
			Offset:     suggestion.Offset,
			Length:     suggestion.Length,
			Snippet:    suggestion.Snippet,
			Reason:     suggestion.Reason,
			Confidence: suggestion.Confidence,
			Repeat:     suggestion.Repeat,
			RepeatRow:  suggestion.RepeatRow,
		})
	}
	return out
}

// DocautoApplySuggestionsRequest names the guesses to write. An empty list
// accepts every suggestion the server still produces.
type DocautoApplySuggestionsRequest struct {
	FieldKeys []string `json:"field_keys"`
}

// --- documents -------------------------------------------------------------

// DocautoDocumentResponse is one processed scan: what was extracted, what is
// wrong with it, what the fill block produced and what the verification block
// found in it.
type DocautoDocumentResponse struct {
	ID            uuid.UUID                 `json:"id"`
	FormVersionID uuid.UUID                 `json:"form_version_id"`
	TaskID        *uuid.UUID                `json:"task_id,omitempty"`
	SourceFileID  *uuid.UUID                `json:"source_file_id,omitempty"`
	OutputFileID  *uuid.UUID                `json:"output_file_id,omitempty"`
	Status        string                    `json:"status"`
	Values        map[string]string         `json:"values"`
	Issues        []docautodom.Issue        `json:"issues"`
	Evidence      map[string]string         `json:"evidence,omitempty"`
	Confidence    map[string]float64        `json:"confidence,omitempty"`
	Disagreements []docautodom.Disagreement `json:"disagreements,omitempty"`
	VerifiedAt    *time.Time                `json:"verified_at,omitempty"`
	ApprovedBy    *uuid.UUID                `json:"approved_by,omitempty"`
	ApprovedAt    *time.Time                `json:"approved_at,omitempty"`
	CreatedAt     time.Time                 `json:"created_at"`
	UpdatedAt     time.Time                 `json:"updated_at"`
}

// DocautoDocumentFromEntity projects a parsed document.
func DocautoDocumentFromEntity(d *docautodom.Document) DocautoDocumentResponse {
	issues := d.Issues
	if issues == nil {
		issues = []docautodom.Issue{}
	}
	values := d.Values
	if values == nil {
		values = map[string]string{}
	}
	disagreements := d.Disagreements
	if disagreements == nil {
		disagreements = []docautodom.Disagreement{}
	}
	return DocautoDocumentResponse{
		ID:            d.ID,
		FormVersionID: d.FormVersionID,
		TaskID:        d.TaskID,
		SourceFileID:  d.SourceFileID,
		OutputFileID:  d.OutputFileID,
		Status:        string(d.Status),
		Values:        values,
		Issues:        issues,
		Evidence:      d.Evidence,
		Confidence:    d.Confidence,
		Disagreements: disagreements,
		VerifiedAt:    d.VerifiedAt,
		ApprovedBy:    d.ApprovedBy,
		ApprovedAt:    d.ApprovedAt,
		CreatedAt:     d.CreatedAt,
		UpdatedAt:     d.UpdatedAt,
	}
}

// UpdateDocautoDocumentRequest corrects extracted values. Only keys of the
// document's form version are accepted.
type UpdateDocautoDocumentRequest struct {
	Values map[string]string `json:"values"`
}

// ApproveDocautoDocumentRequest records the review decision. Reason is
// mandatory when the document still has blocking issues: an override must
// say why.
type ApproveDocautoDocumentRequest struct {
	Reason string `json:"reason"`
}

// --- admin block registry --------------------------------------------------

// AutomationBlockResponse is one row of the superadmin block switch list.
// Kind groups the row in the admin screen (trigger / condition / action); it
// is empty for a stored switch whose type is no longer built in.
type AutomationBlockResponse struct {
	Type      string     `json:"type"`
	Kind      string     `json:"kind,omitempty"`
	Enabled   bool       `json:"enabled"`
	UpdatedBy *uuid.UUID `json:"updated_by,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// AutomationBlockFromEntity projects a registry row. A block that still has
// no row is reported enabled with no audit stamp — that is the default, not
// an edit someone made.
func AutomationBlockFromEntity(b *automationdom.BlockSetting) AutomationBlockResponse {
	resp := AutomationBlockResponse{Type: b.BlockType, Kind: string(b.Kind), Enabled: b.Enabled}
	if !b.UpdatedAt.IsZero() {
		updatedAt := b.UpdatedAt
		resp.UpdatedAt = &updatedAt
		resp.UpdatedBy = b.UpdatedBy
	}
	return resp
}

// UpdateAutomationBlockRequest toggles one block.
type UpdateAutomationBlockRequest struct {
	Enabled bool `json:"enabled"`
}
