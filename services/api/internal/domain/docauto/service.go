package docauto

import (
	"context"

	"github.com/google/uuid"
)

// ParseInput starts a parse run for one task/scan against a form.
// VersionID pins an exact published version; nil means the form's latest
// published version is resolved at run time.
type ParseInput struct {
	ProjectID uuid.UUID
	FormID    uuid.UUID
	VersionID *uuid.UUID
	TaskID    uuid.UUID
	ActorID   uuid.UUID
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

// FormInput creates a draft form. Template is the uploaded docx/xlsx file; it
// is required for docx/xlsx formats and ignored for json.
type FormInput struct {
	Name         string
	Description  string
	OutputFormat OutputFormat
	ParentFormID *uuid.UUID
	Fields       []Field
	Rules        []Rule

	TemplateFileName    string
	TemplateContentType string
	Template            []byte
}

// FormDraftInput updates a draft form. Nil fields stay untouched.
type FormDraftInput struct {
	Name        *string
	Description *string
	Fields      *[]Field
	Rules       *[]Rule

	TemplateFileName    string
	TemplateContentType string
	Template            []byte
	ClearTemplate       bool
}

// Service is the docauto feature's public surface: the HTTP API and the two
// automation blocks both go through it.
type Service interface {
	ListForms(ctx context.Context, projectID uuid.UUID) ([]*Form, error)
	GetForm(ctx context.Context, projectID, formID uuid.UUID) (*Form, error)
	CreateForm(ctx context.Context, projectID, actorID uuid.UUID, in FormInput) (*Form, error)
	UpdateForm(ctx context.Context, projectID, formID, actorID uuid.UUID, in FormDraftInput) (*Form, error)
	PublishForm(ctx context.Context, projectID, formID, actorID uuid.UUID) (*FormVersion, error)

	ParseTaskDocument(ctx context.Context, in ParseInput) (*Document, error)
	FillTaskDocument(ctx context.Context, in FillInput) (*Document, error)
	// FillDocument fills an already parsed document from the review screen;
	// form and task are resolved from the document itself.
	FillDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID) (*Document, error)

	GetDocument(ctx context.Context, projectID, documentID uuid.UUID) (*Document, error)
	// ApproveDocument marks a document reviewed. A document with blocking
	// issues may only be approved with a non-empty overrideReason; the
	// reason is recorded as a warning-level issue so the decision stays
	// auditable on the document itself.
	ApproveDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID, overrideReason string) (*Document, error)
	UpdateDocumentValues(ctx context.Context, projectID, documentID uuid.UUID, values map[string]string) (*Document, error)
}
