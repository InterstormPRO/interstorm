package docauto

import (
	"context"

	"github.com/google/uuid"
)

// Repository is the persistence port for docauto forms, versions and parsed
// documents.
type Repository interface {
	// ListForms returns the project's forms, newest first.
	ListForms(ctx context.Context, projectID uuid.UUID) ([]*Form, error)
	// GetForm loads one form of the project.
	GetForm(ctx context.Context, projectID, formID uuid.UUID) (*Form, error)
	// CreateForm inserts a draft form.
	CreateForm(ctx context.Context, form *Form) error
	// UpdateForm rewrites the editable draft columns.
	UpdateForm(ctx context.Context, form *Form) error
	// PublishForm inserts the next immutable version and marks the form
	// published in one transaction. It fills version.ID and version.Version.
	PublishForm(ctx context.Context, form *Form, version *FormVersion) error
	// GetVersion loads one published version of a form.
	GetVersion(ctx context.Context, formID, versionID uuid.UUID) (*FormVersion, error)
	// GetVersionByID loads a version without knowing its form — a parsed
	// document only stores the version it ran against.
	GetVersionByID(ctx context.Context, versionID uuid.UUID) (*FormVersion, error)
	// LatestVersion returns the newest published version of a form, or
	// ErrNotPublished.
	LatestVersion(ctx context.Context, formID uuid.UUID) (*FormVersion, error)
	// CreateDocument inserts a parsed document.
	CreateDocument(ctx context.Context, doc *Document) error
	// UpdateDocument rewrites values/issues/status/output of a document.
	UpdateDocument(ctx context.Context, doc *Document) error
	// GetDocument loads one document of the project.
	GetDocument(ctx context.Context, projectID, documentID uuid.UUID) (*Document, error)
	// LatestDocumentForTask returns the newest document parsed on a task.
	LatestDocumentForTask(ctx context.Context, projectID, taskID uuid.UUID) (*Document, error)
}
