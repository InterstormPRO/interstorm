package docauto

import (
	"context"

	"github.com/google/uuid"
)

// ParseInput starts a parse run for one task/scan against a form.
// VersionID pins an exact published version; nil means the form's latest
// published version is resolved at run time. Strategy says how fields are
// filled: auto resolves patterns first and asks the model only about the
// rest, rules never calls a model, llm skips the deterministic pass.
type ParseInput struct {
	ProjectID uuid.UUID
	FormID    uuid.UUID
	VersionID *uuid.UUID
	TaskID    uuid.UUID
	ActorID   uuid.UUID
	Strategy  ExtractionStrategy
}

// FillInput starts a fill run for a parsed document (DocumentID nil = the
// newest document parsed on the task).
type FillInput struct {
	ProjectID  uuid.UUID
	FormID     uuid.UUID
	TaskID     uuid.UUID
	ActorID    uuid.UUID
	DocumentID *uuid.UUID
}

// VerifyInput starts a verification run: the document (nil = the newest one on
// the task) is compared with its form's values, the scan it was parsed from and
// the file the fill block produced. FormID is only used for the block's own
// bookkeeping; the checks read the form version the document was parsed
// against.
type VerifyInput struct {
	ProjectID  uuid.UUID
	FormID     *uuid.UUID
	TaskID     uuid.UUID
	ActorID    uuid.UUID
	DocumentID *uuid.UUID
}

// FormInput creates a draft form. Template is the uploaded docx/xlsx file; it
// is required for docx/xlsx formats and ignored for json. JSONTemplate is the
// uploaded JSON structure a json form's output repeats, so the two are
// alternatives chosen by OutputFormat.
type FormInput struct {
	Name              string
	Description       string
	OutputFormat      OutputFormat
	ParentFormID      *uuid.UUID
	Fields            []Field
	Repeats           []Repeat
	Rules             []Rule
	CoverageThreshold int

	TemplateFileName    string
	TemplateContentType string
	Template            []byte

	JSONTemplate []byte
}

// FormDraftInput updates a draft form. Nil fields stay untouched.
type FormDraftInput struct {
	Name              *string
	Description       *string
	Fields            *[]Field
	Repeats           *[]Repeat
	Rules             *[]Rule
	CoverageThreshold *int

	TemplateFileName    string
	TemplateContentType string
	Template            []byte
	ClearTemplate       bool

	// JSONTemplate replaces a json form's structure; ClearJSONTemplate drops
	// it, which makes the filler fall back to a flat key → value object.
	JSONTemplate      []byte
	ClearJSONTemplate bool
}

// Service is the docauto feature's public surface: the HTTP API and the two
// automation blocks both go through it.
type Service interface {
	ListForms(ctx context.Context, projectID uuid.UUID) ([]*Form, error)
	GetForm(ctx context.Context, projectID, formID uuid.UUID) (*Form, error)
	CreateForm(ctx context.Context, projectID, actorID uuid.UUID, in FormInput) (*Form, error)
	UpdateForm(ctx context.Context, projectID, formID, actorID uuid.UUID, in FormDraftInput) (*Form, error)
	// PublishForm freezes the draft as the next version. The returned missing
	// tokens are the fields' placeholders the template does not contain — the
	// version is still published (a placeholder may be added to the template
	// later), but the editor warns that those values would not be written.
	PublishForm(ctx context.Context, projectID, formID, actorID uuid.UUID) (*FormVersion, []string, error)

	ParseTaskDocument(ctx context.Context, in ParseInput) (*Document, error)
	FillTaskDocument(ctx context.Context, in FillInput) (*Document, error)
	// VerifyTaskDocument checks a filled document against the scan it was
	// parsed from and the file the fill produced, stores the disagreements
	// on the document and attaches the протокол разногласий to the task when
	// there are any.
	VerifyTaskDocument(ctx context.Context, in VerifyInput) (*Document, error)
	// FillDocument fills an already parsed document from the review screen;
	// form and task are resolved from the document itself.
	FillDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID) (*Document, error)
	// VerifyDocument re-runs the check from the review screen, on a document
	// the fill block already produced.
	VerifyDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID) (*Document, error)

	GetDocument(ctx context.Context, projectID, documentID uuid.UUID) (*Document, error)
	// LatestTaskDocument returns the newest document the blocks produced on
	// the task (ErrDocumentNotFound when there is none). The automation engine
	// reads it back after a block ran to publish {{docauto.*}} template vars —
	// see worker.automationDocautoRunner.
	LatestTaskDocument(ctx context.Context, projectID, taskID uuid.UUID) (*Document, error)
	// DocumentOutputFile returns the file the fill block produced for a
	// document — its bytes, the name it was attached under and its content
	// type — so the send block can put the file itself on the wire. A document
	// that has not been filled yet is ErrNotFilled.
	DocumentOutputFile(ctx context.Context, projectID, documentID uuid.UUID) (fileName, contentType string, data []byte, err error)
	// TaskDocument resolves the document a block works on: the pinned one when
	// documentID is set, otherwise the newest the blocks produced on the task
	// (ErrDocumentNotFound when there is none). A pinned document that belongs
	// to another task is ErrInvalidInput, so a node can never hand on a
	// document from a task it was not pointed at.
	TaskDocument(ctx context.Context, projectID, taskID uuid.UUID, documentID *uuid.UUID) (*Document, error)
	// ApproveDocument marks a document reviewed. A document with blocking
	// issues may only be approved with a non-empty overrideReason; the
	// reason is recorded as a warning-level issue so the decision stays
	// auditable on the document itself.
	ApproveDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID, overrideReason string) (*Document, error)
	UpdateDocumentValues(ctx context.Context, projectID, documentID uuid.UUID, values map[string]string) (*Document, error)

	// GetFormMarkup returns the template's blocks — in body order, with the
	// tokens already in it and, when the preview could be rendered, the box
	// each block occupies on the page. It is the Studio editor's read.
	GetFormMarkup(ctx context.Context, projectID, formID uuid.UUID) (*MarkupMap, error)
	// FormMarkupPreview renders the template to PDF for the editor's canvas.
	// ErrProviderNotConfigured means office conversion is unavailable: the
	// editor then shows the structure tree only.
	FormMarkupPreview(ctx context.Context, projectID, formID uuid.UUID) (*MarkupPreview, error)
	// MarkFormField writes a field's placeholder over a selection of a block.
	// ErrMarkupStale means the block or the field is gone.
	MarkFormField(ctx context.Context, projectID, formID, actorID uuid.UUID, edit MarkupTokenEdit) (*Form, error)
	// UnmarkFormField removes a field's placeholder from the template.
	UnmarkFormField(ctx context.Context, projectID, formID, actorID uuid.UUID, fieldKey string) (*Form, error)
	// RebindFormField moves a field's placeholder: the old one is removed and a
	// new one is written at the given position.
	RebindFormField(ctx context.Context, projectID, formID, actorID uuid.UUID, edit MarkupTokenEdit) (*Form, error)
	// MarkFormRepeat turns a template row into a repeating group.
	MarkFormRepeat(ctx context.Context, projectID, formID, actorID uuid.UUID, edit MarkupRepeatEdit) (*Form, error)
	// UnmarkFormRepeat removes a group's markers from the template.
	UnmarkFormRepeat(ctx context.Context, projectID, formID, actorID uuid.UUID, group string) (*Form, error)
	// BindFormFieldPath points a field at a path of the JSON template, which is
	// how a json form is marked up instead of tokens.
	BindFormFieldPath(ctx context.Context, projectID, formID, actorID uuid.UUID, binding MarkupJSONBinding) (*Form, error)
	// ResetFormMarkup restores the template from the original upload, dropping
	// every token and repeat marker the editor wrote.
	ResetFormMarkup(ctx context.Context, projectID, formID, actorID uuid.UUID) (*Form, error)
	// SuggestFormMarkup reports the places the system can work out for itself
	// from the template's own text and the field definitions: it is the preview
	// the editor shows before anything is written, and it writes nothing.
	SuggestFormMarkup(ctx context.Context, projectID, formID uuid.UUID) (*MarkupSuggestions, error)
	// ApplyMarkupSuggestions writes the accepted suggestions in one pass over
	// the template. fieldKeys selects them by field key; empty accepts all.
	ApplyMarkupSuggestions(ctx context.Context, projectID, formID, actorID uuid.UUID, fieldKeys []string) (*Form, error)
}
